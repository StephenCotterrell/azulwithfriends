import assert from 'node:assert/strict';
import test from 'node:test';
import { planOpponentDraft } from '../../web/src/opponentDraft.ts';

const factory = (index) => ({ kind: 'factory', source: 1, index });
const floor = (index) => ({ kind: 'floor', index });
const center = (color) => ({ kind: 'center', color });
const pattern = (row, index) => ({ kind: 'pattern', row, index });

function positions({ source = 1, color = 'blue', row = 1, count = 2, variant = 5 } = {}) {
  const move = { source, color, row };
  const before = {
    matchId: 'room:1', revision: 4, round: 1, turn: 2, finished: false, variant,
    factories: [['red', 'blue', 'black', 'blue'], ...Array.from({ length: variant - 1 }, () => [])],
    center: ['yellow'], markerInCenter: true,
    legalMoves: [move], players: [{}, { floor: [], lines: Array.from({ length: variant }, () => ({ color: '', count: 0 })) }],
  };
  const after = structuredClone(before);
  Object.assign(after, { lastMove: { ...move, count, seat: 2 }, revision: 5, turn: 1 });
  return { before, after };
}

test('a factory draft fills the row, spills excess to the floor and moves leftovers to the center', () => {
  const { before, after } = positions();
  after.factories[0] = [];
  after.center = ['yellow', 'red', 'black'];
  after.players[1].lines[0] = { color: 'blue', count: 1 };
  after.players[1].floor = ['blue'];
  assert.deepEqual(planOpponentDraft(before, after, 1), [
    { tile: 'red', from: factory(0), to: center('red') },
    { tile: 'blue', from: factory(1), to: pattern(1, 0) },
    { tile: 'black', from: factory(2), to: center('black') },
    { tile: 'blue', from: factory(3), to: floor(0) },
  ]);

  for (const change of [{ revision: 6 }, { round: 2 }, { matchId: 'room:9' }, { finished: true }, { turn: 2 }, { lastMove: null }]) {
    assert.deepEqual(planOpponentDraft(before, { ...after, ...change }, 1), []);
  }
  assert.deepEqual(planOpponentDraft(before, after, 2), []);
  assert.deepEqual(planOpponentDraft(before, { ...after, center: [] }, 1), []);
});

test('the first center draft claims the marker before overflow and never invents a floor slot', () => {
  const { before, after } = positions({ source: 0, color: 'purple', row: 7, count: 3, variant: 7 });
  before.center = ['purple', 'yellow', 'purple', 'purple'];
  before.players[1].lines[6] = { color: 'purple', count: 6 };
  before.players[1].floor = Array(5).fill('green');
  after.center = ['yellow'];
  after.markerInCenter = false;
  after.players[1].lines[6] = { color: 'purple', count: 7 };
  after.players[1].floor = [...before.players[1].floor, 'first', 'purple'];

  const draft = planOpponentDraft(before, after, 1);
  assert.deepEqual(draft, [
    { tile: 'first', from: { kind: 'centerMarker' }, to: floor(5) },
    { tile: 'purple', from: center('purple'), to: pattern(7, 0) },
    { tile: 'purple', from: center('purple'), to: floor(6) },
    { tile: 'purple', from: center('purple'), to: { kind: 'discard' } },
  ]);

  before.players[1].floor = after.players[1].floor = Array(7).fill('green');
  const fullFloor = planOpponentDraft(before, after, 1);
  assert.deepEqual(fullFloor.map(({ to }) => to.kind), ['freeMarker', 'pattern', 'discard', 'discard']);
});
