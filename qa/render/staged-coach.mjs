// The signed Labs browser harness supplies a real shuffled room and a local
// explanation provider. Gameplay and authorization always use the production API.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';

const panel = page => page.getByRole('region', {name: 'Tentative draft'});
const mode = page => page.getByRole('switch', {name: 'Coach mode'});
const keep = page => panel(page).getByRole('button', {name: 'Keep move', exact: true});
const more = page => panel(page).getByRole('button', {name: 'Explain with AI', exact: true});
const pathOf = request => new URL(request.url()).pathname;
const until = (page, path) => page.waitForResponse(r => pathOf(r) === path && r.request().method() === 'POST');
const atRevision = (page, revision) => page.locator(`.game-table[data-game-revision="${revision}"]`);

async function json(response) {
  assert.equal(response.status(), 200, `${pathOf(response)} returned ${response.status()}`);
  return response.json();
}

async function snapshot(page, path) {
  const [room, history] = await Promise.all([path, path + '/history'].map(async p => json(await page.request.get(p))));
  return {room, history};
}

async function activate(page, button, keyboard) {
  if (keyboard) {
    await button.focus();
    await page.keyboard.press('Enter');
  } else await button.tap();
}

async function stage(page, path, game, move, keyboard) {
  const group = page.locator(`button.tile-group[data-source="${move.source}"][data-color="${move.color}"]:enabled`).first();
  if (await group.getAttribute('aria-pressed') !== 'true') await activate(page, group, keyboard);
  const response = until(page, path);
  const scrollAtPlacement = page.evaluate(() => new Promise(done =>
    document.addEventListener('click', () => done(window.scrollY), {once: true, capture: true})));
  await activate(page, page.locator(`.own button[data-row="${move.row}"]:enabled`), keyboard);
  const reply = await response;
  assert.deepEqual(reply.request().postDataJSON(), {matchId: game.matchId, revision: game.revision, move});
  const advice = await json(reply);
  assert.equal(advice.matchId, game.matchId);
  assert.equal(advice.revision, game.revision);
  assert.equal(advice.round, game.round);
  assert.equal(advice.explanationAvailable, true);
  assert(advice.receipt);
  assert.deepEqual(advice.played.branch.move, move);
  assert.deepEqual(advice.played.preview.move, move);
  if (advice.alternative) {
    const alt = advice.alternative.branch.move;
    assert.notDeepEqual(alt, move);
    assert(game.legalMoves.some(legal => legal.source === alt.source && legal.color === alt.color && legal.row === alt.row));
  }
  assert(!Object.keys(advice).some(key => /reply|bag|refill/i.test(key)), 'stage revealed an opponent reply or hidden supply');
  const supply = advice.played.supply;
  const rest = game.factories[move.source - 1].filter(color => color !== move.color);
  assert.deepEqual(supply.factories, game.factories.map((tiles, i) => i === move.source - 1 ? [] : tiles));
  assert.deepEqual(supply.center, [...game.center, ...rest]);
  assert.equal(supply.markerInCenter, game.markerInCenter);
  await panel(page).waitFor();
  if (keyboard) {
    assert(await panel(page).getByRole('heading', {name: 'Tentative draft'}).evaluate(el => el === document.activeElement), 'a keyboard stage lost review focus');
  }
  const board = page.locator('[data-staged-board]');
  await board.waitFor();
  assert(await keep(page).isEnabled(), 'engine review did not enable Keep');
  assert.equal(await page.locator('[data-live-bot-result], [data-live-coach-report]').count(), 0);
  const palette = ['blue', 'yellow', 'red', 'black', 'white', 'first'];
  const readTiles = tiles => tiles.evaluateAll((nodes, colors) => nodes.map(n => colors.find(c => n.classList.contains(c)) || ''), palette);
  const preview = advice.played.preview;
  for (const [i, line] of preview.lines.entries()) {
    const slots = board.locator(`[data-row="${i + 1}"] .pattern-tiles .ceramic`);
    const expected = Array(i + 1 - line.count).fill('').concat(Array(line.count).fill(line.color));
    assert.deepEqual(await readTiles(slots), expected, 'the normal human board did not render its tentative line');
  }
  const floor = await readTiles(board.locator('.floor li .ceramic'));
  assert.deepEqual(floor, preview.floor.concat(Array(7 - preview.floor.length).fill('')));
  const wall = await board.locator('.wall-row .ceramic').evaluateAll(cells => cells.map(cell => !cell.classList.contains('ghost')));
  assert.deepEqual(wall, game.players[0].wall.flat(), 'the tentative board prematurely scored its wall');
  assert.equal(await board.locator('.ceramic[data-preview-arrival]').count(),
    advice.played.branch.placed + advice.played.branch.toFloor + Number(advice.played.branch.markerToFloor));
  const rack = page.getByRole('region', {name: 'Drafting area'});
  for (const [i, factory] of supply.factories.entries()) {
    const tiles = rack.locator(`.factory-rack button[data-source="${i + 1}"]`);
    assert.deepEqual(await tiles.evaluateAll(nodes => nodes.map(n => n.dataset.color)), factory);
  }
  const centers = await rack.locator('.center-groups button').evaluateAll(nodes => nodes.map(node => node.getAttribute('aria-label')));
  const expectedCenter = palette.filter(c => supply.center.includes(c))
    .map(c => `Take ${supply.center.filter(tile => tile === c).length} ${c} from Center`);
  assert.deepEqual(centers, expectedCenter, 'visible center differs from the after-placement supply');
  assert.equal(await rack.locator('button.tile-group:enabled').count(), 0);
  const lesson = advice.facts.find(f => f.id === 'comparison') ?? advice.facts.find(f => f.id === 'played.score');
  assert((await panel(page).innerText()).includes(lesson.text), 'the rule-based coaching did not match the grounded engine fact');
  return {advice, scroll: await scrollAtPlacement};
}

async function tryAgain(page, move, keyboard, scroll) {
  await activate(page, panel(page).getByRole('button', {name: 'Try again', exact: true}), keyboard);
  await panel(page).waitFor({state: 'hidden'});
  assert.equal(await page.locator('[data-staged-board]').count(), 0);
  const destination = page.locator(`.own button[data-row="${move.row}"]:enabled`);
  assert(await destination.evaluate(el => el === document.activeElement), 'Try again lost the original destination focus');
  assert(Math.abs(await page.evaluate(() => window.scrollY) - scroll) <= 1, 'Try again lost the original board scroll position');
  assert.equal(await page.locator(`.tile-group[data-source="${move.source}"][data-color="${move.color}"]`).first().getAttribute('aria-pressed'), 'true');
}

async function screenshot(page, width) {
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
  const dir = process.env.AZUL_STAGED_COACH_SCREENSHOTS;
  if (!dir) return;
  await mkdir(dir, {recursive: true});
  await page.screenshot({path: join(dir, `staged-coach-${width}.png`), fullPage: true});
}

async function deny(page, path, data, headers, code) {
  for (const action of ['', '/explain', '/keep']) {
    const body = {...data};
    if (!action) delete body.receipt;
    const denied = await page.request.post(path + action, {headers, data: body});
    assert.equal(denied.status(), code, `authorization on ${path + action}`);
    assert(!Object.hasOwn(await denied.json(), 'played'));
  }
}

export async function checkStageOwner(page, room, owner, otherOwner) {
  const game = (await json(await page.request.get('/api/rooms/' + room.id))).game;
  const base = '/api/labs/rooms/' + room.id + '/coach/stage';
  const body = {matchId: game.matchId, revision: game.revision, move: game.legalMoves[0]};
  const report = await json(await page.request.post(base, {data: body, headers: {Authorization: 'Bearer ' + owner.token}}));
  assert.equal(report.explanationAvailable, false, 'the ordinary deterministic fixture should be usable with AI disabled');
  await deny(page, base, {...body, receipt: report.receipt}, {Authorization: 'Bearer ' + otherOwner.token}, 404);
}

export async function checkStagedCoach(page, start, owner, denied) {
  await page.setViewportSize({width: 1280, height: 900});
  const posts = [];
  page.on('request', r => { if (r.method() === 'POST') posts.push(pathOf(r)); });
  const room = await start(page);
  const path = '/api/rooms/' + room.id;
  const base = '/api/labs/rooms/' + room.id + '/coach/stage';
  const before = await snapshot(page, path);
  const game = before.room.game;
  const toggle = mode(page);
  await toggle.waitFor();
  assert.equal(await toggle.getAttribute('aria-checked'), 'false');
  await activate(page, toggle, true);
  assert.equal(await toggle.getAttribute('aria-checked'), 'true');
  const candidates = game.legalMoves.filter(m => m.row === 1 && m.source > 0);
  const take = m => game.factories[m.source - 1].filter(c => c === m.color).length;
  const second = candidates.reduce((best, m) => take(m) > take(best) ? m : best);
  const first = {...second, row: 2};
  const final = {...first, row: 0};
  const opponent = page.locator('.opponent-overview [data-draft-seat="2"]');
  const opponentTiles = () => opponent.locator('.ceramic').evaluateAll(tiles => tiles.map(tile => tile.className));
  const originalOpponent = await opponentTiles();
  assert(originalOpponent.length > 0);
  const {advice: firstReport, scroll: desktopScroll} = await stage(page, base, game, first, true);
  assert.deepEqual(await opponentTiles(), originalOpponent, 'stage altered the opponent’s board');
  assert.equal(posts.filter(p => p === base + '/explain').length, 0, 'a stage dispatched an implicit model request');
  await screenshot(page, 1280);
  const signedRequest = {matchId: game.matchId, revision: game.revision, move: first, receipt: firstReport.receipt};
  await deny(page, base, signedRequest, {}, 401);
  await deny(page, base, signedRequest, {Authorization: 'Bearer ' + denied.token}, 403);
  const foreign = await page.context().browser().newContext({baseURL: new URL(page.url()).origin});
  try {
    const visitor = await foreign.newPage();
    assert.equal((await visitor.request.post('/api/session/guest', {data: {}})).status(), 201);
    await deny(visitor, base, signedRequest, {Authorization: 'Bearer ' + owner.token}, 403);
  } finally { await foreign.close(); }

  // The fake provider fails this explicit request. The rule-based review and
  // both decision controls must remain usable.
  const failed = until(page, base + '/explain');
  await activate(page, more(page), true);
  const failure = await failed;
  assert(failure.status() >= 500, 'expected the local provider failure to be reported');
  await panel(page).locator('[data-stage-explain-status]').filter({hasText: /unavailable/i}).waitFor();
  assert(await keep(page).isEnabled());
  await tryAgain(page, first, true, desktopScroll);
  assert.deepEqual(await snapshot(page, path), before, 'Try again changed the room, draw state visible to players, or replay');

  // Deliver a genuine authorized fake-provider result only after a different
  // move is being reviewed at the very same match and board revision.
  await page.setViewportSize({width: 390, height: 844});
  const {advice: secondReport, scroll: mobileScroll} = await stage(page, base, game, second, false);
  const rect = async locator => {
    const box = await locator.boundingBox();
    return [Math.round(box.y), Math.round(box.y + box.height)].join('–');
  };
  console.log('390px touch, line 1 before action scrolling: board y=' + await rect(page.locator('[data-staged-board]')) +
    ', review y=' + await rect(panel(page)) + ', decision buttons y=' + await rect(panel(page).locator('.stage-actions')) + ', viewport height 844.');
  const actions = await panel(page).locator('.stage-actions').boundingBox();
  assert(actions.y >= -1 && actions.y + actions.height <= 845, 'mobile stage actions were outside the visible viewport');
  const ready = Promise.withResolvers(), release = Promise.withResolvers(), delivered = Promise.withResolvers();
  await page.route(url => url.pathname === base + '/explain', async route => {
    try {
      const response = await route.fetch();
      assert.deepEqual((await json(response)).move, second);
      ready.resolve();
      await release.promise;
      await route.fulfill({response});
      delivered.resolve();
    } catch (error) { ready.reject(error); delivered.resolve(error); }
  }, {times: 1});
  let finalReport;
  try {
    await more(page).click();
    await ready.promise;
    assert(await keep(page).isEnabled(), 'a pending optional explanation blocked Keep');
    await tryAgain(page, second, false, mobileScroll);
    ({advice: finalReport} = await stage(page, base, game, final, false));
    assert.notEqual(finalReport.receipt, secondReport.receipt);
    release.resolve();
    const error = await delivered.promise;
    if (error) throw error;
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.equal(await panel(page).locator('[data-stage-explanation]').count(), 0, 'old explanation leaked into the new move');
  } finally { release.resolve(); }

  const explained = until(page, base + '/explain');
  await more(page).click();
  const answer = await json(await explained);
  assert.deepEqual(answer.move, final);
  const grounded = finalReport.facts.find(f => f.id === 'played.score').text;
  assert.deepEqual(answer.statements, [grounded]);
  await panel(page).locator('[data-stage-explanation]').getByText(grounded, {exact: true}).waitFor();
  await screenshot(page, 390);
  assert.deepEqual(await snapshot(page, path), before, 'stage or explanation advanced the revision or the bot');
  assert.deepEqual(await opponentTiles(), originalOpponent);
  assert(!posts.some(p => p.endsWith('/moves') || p.endsWith('/bot-pick') || p.endsWith('/coach')));
  assert.equal(posts.filter(p => p === base + '/keep').length, 0);

  // Hold the real commit response across a double click. The history is the
  // final authority on how many drafts were committed.
  const commit = until(page, base + '/keep');
  const releaseCommit = Promise.withResolvers();
  await page.route(url => url.pathname === base + '/keep', async route => {
    const response = await route.fetch();
    await releaseCommit.promise;
    await route.fulfill({response});
  }, {times: 1});
  try {
    await keep(page).dblclick();
  } finally { releaseCommit.resolve(); }
  const response = await commit;
  assert.deepEqual(response.request().postDataJSON(), {matchId: game.matchId, revision: game.revision, move: final, receipt: finalReport.receipt});
  const saved = await json(response);
  await atRevision(page, saved.game.revision).waitFor();
  await panel(page).waitFor({state: 'hidden'});
  const after = await snapshot(page, path);
  const drafts = after.history.events.slice(before.history.events.length).filter(e => e.kind === 'draft').map(e => e.table.lastMove);
  assert.deepEqual(drafts.map(move => move.seat), [1, 2]);
  assert.equal(drafts[0].source, final.source);
  assert.equal(drafts[0].color, final.color);
  assert.equal(drafts[0].row, final.row);
  assert.equal(posts.filter(p => p === base + '/keep').length, 1);
  assert(!posts.some(p => p.endsWith('/moves')), 'staged review also submitted a public move');
  assert.equal(posts.filter(p => p === base + '/explain').length, 3);
  const undo = page.waitForResponse(r => pathOf(r).endsWith('/undo') && r.request().method() === 'POST');
  await page.getByRole('button', {name: 'Undo', exact: true}).click();
  const restored = await json(await undo);
  await atRevision(page, restored.game.revision).waitFor();
  for (const key of ['matchId', 'round', 'turn', 'players', 'factories', 'center', 'markerInCenter', 'lastMove']) {
    assert.deepEqual(restored.game[key], game[key], 'Undo failed to restore ' + key);
  }
  assert.equal(restored.game.canUndo, false);
  assert.deepEqual((await snapshot(page, path)).history.events, before.history.events);
  console.log('Staged practice: keyboard + 390px board, three explicit local explanations, stale result isolation, one protected Keep and bot reply, exact Try again and Undo restoration.');
}
