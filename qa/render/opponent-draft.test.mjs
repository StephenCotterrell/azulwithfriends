import assert from 'node:assert/strict';
import test from 'node:test';
import { planDraft, planOpponentDraft } from '../../web/src/opponentDraft.ts';

const factory = (index) => ({ kind: 'factory', source: 1, index });
const floor = (index, seat = 2) => ({ kind: 'floor', seat, index });
const center = (color) => ({ kind: 'center', color });
const pattern = (row, index, seat = 2) => ({ kind: 'pattern', seat, row, index });

function positions({ source = 1, color = 'blue', row = 1, count = 2, variant = 5, seat = 2 } = {}) {
  const move = { source, color, row };
  const board = () => ({
    score: 0, bonus: { rows: 0, columns: 0, colors: 0 }, floor: [],
    lines: Array.from({ length: variant }, () => ({ color: '', count: 0 })),
    wall: Array.from({ length: variant }, () => Array(variant).fill(false)),
  });
  const before = {
    matchId: 'room:1', revision: 4, round: 1, turn: seat, finished: false, variant, winners: [],
    factories: [['red', 'blue', 'black', 'blue'], ...Array.from({ length: variant - 1 }, () => [])],
    center: ['yellow'], markerInCenter: true,
    legalMoves: [move], players: [board(), board()],
  };
  const after = structuredClone(before);
  Object.assign(after, { lastMove: { ...move, count, seat }, revision: 5, turn: 3 - seat });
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

  const unrelatedBoardChange = structuredClone(after);
  unrelatedBoardChange.players[0].floor.push('yellow');
  assert.deepEqual(planDraft(before, unrelatedBoardChange), []);

  const unrelatedLineChange = structuredClone(after);
  unrelatedLineChange.players[1].lines[1] = { color: 'red', count: 1 };
  assert.deepEqual(planDraft(before, unrelatedLineChange), []);

  const scored = structuredClone(after);
  scored.players[1].wall[1][0] = true;
  assert.deepEqual(planDraft(before, scored), []);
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
    { tile: 'purple', from: center('purple'), to: { kind: 'discard', seat: 2 } },
  ]);

  before.players[1].floor = after.players[1].floor = Array(7).fill('green');
  const fullFloor = planOpponentDraft(before, after, 1);
  assert.deepEqual(fullFloor.map(({ to }) => to.kind), ['freeMarker', 'pattern', 'discard', 'discard']);
});

test('a confirmed player draft can supply the center tiles and marker for a consecutive confirmed bot draft', () => {
  const { before, after: intermediate } = positions({ color: 'red', count: 1, seat: 1 });
  delete intermediate.legalMoves;
  intermediate.factories[0] = [];
  intermediate.center = ['yellow', 'blue', 'black', 'blue'];
  intermediate.players[0].lines[0] = { color: 'red', count: 1 };
  const after = structuredClone(intermediate);
  Object.assign(after, {
    revision: 6, turn: 1, markerInCenter: false, center: ['yellow', 'black'],
    lastMove: { source: 0, color: 'blue', row: 1, seat: 2, count: 2 },
  });
  after.players[1].lines[0] = { color: 'blue', count: 1 };
  after.players[1].floor = ['first', 'blue'];

  assert.deepEqual(planDraft(before, intermediate), [
    { tile: 'red', from: factory(0), to: pattern(1, 0, 1) },
    { tile: 'blue', from: factory(1), to: center('blue') },
    { tile: 'black', from: factory(2), to: center('black') },
    { tile: 'blue', from: factory(3), to: center('blue') },
  ]);
  assert.deepEqual(planDraft(intermediate, after), [
    { tile: 'first', from: { kind: 'centerMarker' }, to: floor(0) },
    { tile: 'blue', from: center('blue'), to: pattern(1, 0) },
    { tile: 'blue', from: center('blue'), to: floor(1) },
  ]);
  assert.deepEqual(planDraft(before, after), [], 'the final reply alone does not prove either adjacent draft');
  assert.deepEqual(planOpponentDraft(before, intermediate, 1), []);
  assert.deepEqual(planOpponentDraft(intermediate, after, 1), planDraft(intermediate, after));
});

test('an unscored history snapshot that exhausts the offers is a round boundary', () => {
  const { before, after } = positions({ source: 0, color: 'yellow', row: 0, count: 1, seat: 1 });
  before.factories[0] = [];
  after.factories[0] = [];
  after.players[0].floor = ['first', 'yellow'];
  after.center = [];
  after.markerInCenter = false;
  assert.deepEqual(planDraft(before, after), []);
});
