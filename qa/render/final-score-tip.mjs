// Production results and immutable archives, via the signed Labs browser harness.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';

const card = page => page.getByRole('region', {name: 'Coach tip', exact: true});
const pathOf = value => decodeURIComponent(new URL(value).pathname);
const tipPath = id => '/api/labs/matches/' + id + '/final-score-tip';
const untilTip = (page, id) => page.waitForResponse(r => pathOf(r.url()) === tipPath(id));

async function capture(page, view) {
  const dir = process.env.AZUL_FINAL_TIP_SCREENSHOTS;
  if (!dir) return;
  await mkdir(dir, {recursive: true});
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.screenshot({path: join(dir, `final-score-tip-${view}.png`), fullPage: true});
}

async function inspectTip(page, history, receipt, width) {
  assert.equal(receipt.matchId, history.matchId);
  assert.equal(receipt.revision, history.revision);
  const {tip} = receipt;
  const before = history.events[tip.preEventIndex];
  const played = history.events[tip.draftEventIndex];
  assert.equal(tip.preEventIndex + 1, tip.draftEventIndex);
  assert.equal(before.table.turn, 1);
  assert.equal(before.table.round, tip.round);
  assert.equal(played.kind, 'draft');
  const {source, color, row, count, seat} = played.table.lastMove;
  assert.equal(seat, 1);
  assert.deepEqual(tip.actual.move, {source, color, row});
  assert.equal(tip.actual.taken, count);
  assert.notDeepEqual(tip.actual.move, tip.alternative.move);

  const panel = card(page);
  await panel.waitFor();
  assert.equal(await panel.count(), 1);
  await panel.getByText(tip.reason, {exact: true}).waitFor();
  for (const [kind, label] of [['actual', 'Your move'], ['alternative', 'Try instead']]) {
    const branch = tip[kind];
    const from = branch.move.source ? 'factory ' + branch.move.source : 'center';
    const to = branch.move.row ? 'line ' + branch.move.row : 'floor';
    const text = (await panel.locator(`[data-tip-branch="${kind}"]`).innerText()).toLowerCase();
    for (const value of [label.toLowerCase(), from, to, branch.move.color, String(branch.taken)]) {
      assert(text.includes(value), 'the displayed move differs from the response: ' + text);
    }
  }
  const scoreText = await panel.locator('[data-tip-scores]').innerText();
  assert.match(scoreText, tip.horizon === 'round-end' ? /round.end/i : /before endgame bonuses/i);
  const shown = scoreText.match(/\d+/g).map(Number);
  assert(shown.includes(tip.actual.score) && shown.includes(tip.alternative.score));
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, 'result overflowed the viewport');
  await capture(page, width === 1280 ? 'room-1280' : width);

  const open = panel.getByRole('button', {name: 'See this turn'});
  await open.focus();
  const scrollBeforeReplay = await page.evaluate(() => window.scrollY);
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', {name: 'Match replay'});
  const board = dialog.locator('[data-history-board]');
  await board.waitFor();
  assert.equal(await board.getAttribute('data-history-index'), String(tip.preEventIndex));
  assert.equal(await board.getAttribute('data-history-kind'), before.kind);
  assert.equal(await board.locator('[data-replay-seat="1"]').getAttribute('aria-pressed'), 'true');
  const human = before.table.players[0];
  const colors = ['blue', 'yellow', 'red', 'black', 'white'];
  const savedWall = human.wall.flatMap((line, r) => line.map((filled, c) =>
    `Wall row ${r + 1}, ${colors[(c - r + 5) % 5]}, ${filled ? 'filled' : 'empty'}`));
  const wall = await board.locator('.history-wall [role=img]').evaluateAll(cells =>
    cells.map(cell => cell.getAttribute('aria-label').split(', added')[0]));
  assert.deepEqual(wall, savedWall, 'the displayed wall must be the human board before this archived draft');
  assert(await board.locator('.history-supply').evaluate(details => details.open));
  await dialog.getByRole('button', {name: 'Next', exact: true}).focus();
  await page.keyboard.press('Enter');
  await dialog.locator(`[data-history-index="${tip.draftEventIndex}"][data-history-kind="draft"]`).waitFor();
  await dialog.getByRole('heading', {name: new RegExp(`took ${count} ${color}$`)}).waitFor();
  if (width === 390) {
    await dialog.getByRole('button', {name: 'Final scores'}).focus();
    await page.keyboard.press('Enter');
  } else await page.keyboard.press('Escape');
  await dialog.waitFor({state: 'detached'});
  assert(await open.evaluate(button => button === document.activeElement), 'anchored replay lost keyboard focus');
  const returnedScroll = await page.evaluate(() => window.scrollY);
  assert(Math.abs(returnedScroll - scrollBeforeReplay) <= 1, 'closing the replay lost the reader’s place');
  console.log(`${width}px tip in round ${tip.round}: archived events ${tip.preEventIndex} → ${tip.draftEventIndex}; ${tip.horizon} totals ${tip.actual.score}/${tip.alternative.score}; focus restored, scroll ${scrollBeforeReplay} → ${returnedScroll}.`);
}

export async function checkFinalScoreTip(page, room, match, {identity, otherInvitee}) {
  const {history, roomURL, path} = match;
  const id = history.matchId;
  const encoded = encodeURIComponent(id);
  const route = '/api/labs/matches/' + encoded + '/final-score-tip';
  const sessionCookie = {name: '__session', value: identity.token, url: new URL(page.url()).origin + '/', sameSite: 'Lax'};
  await page.context().addCookies([sessionCookie]);
  await page.setViewportSize({width: 1280, height: 900});
  const firstRead = untilTip(page, id);
  await page.goto(roomURL);
  const initial = await firstRead;
  assert.equal(initial.status(), 200);
  assert((await initial.request().headerValue('authorization')) === 'Bearer ' + identity.token);
  assert.match(initial.headers()['cache-control'], /no-store/);
  const receipt = await initial.json();
  await inspectTip(page, history, receipt, 1280);
  const fresh = await page.request.get(path + '/history');
  assert.deepEqual(await fresh.json(), history, 'using the tip wrote to the replay');
  assert.equal((await page.request.get(route)).status(), 401, 'guest cookies alone opened the private tip');
  const foreign = await page.request.get(route, {headers: {Authorization: 'Bearer ' + otherInvitee.token}});
  assert.equal(foreign.status(), 404, 'a second invited identity used the owner’s browser history');
  assert(!Object.hasOwn(await foreign.json(), 'tip'));

  // Simulate a browser that lost its local storage. Archived ownership must
  // remain authoritative, and signed-out results must still avoid tip reads.
  const browserArchive = '/my-games/' + encoded + '/results';
  await page.context().clearCookies({name: '__session'});
  await page.evaluate(() => localStorage.clear());
  const browserCalls = [];
  const watchBrowser = request => {
    const path = pathOf(request.url());
    if (path.startsWith('/api/labs') || path.includes('/Clerk')) browserCalls.push(path);
  };
  page.on('request', watchBrowser);
  await page.goto(browserArchive);
  await page.getByRole('region', {name: 'Game result'}).waitFor();
  assert.equal(await card(page).count(), 0);
  assert.deepEqual(browserCalls, []);
  page.off('request', watchBrowser);
  await page.context().addCookies([sessionCookie]);
  const remembered = untilTip(page, id);
  await page.reload();
  const saved = await remembered;
  assert.equal(saved.status(), 200);
  assert.deepEqual(await saved.json(), receipt);
  await card(page).waitFor();
  assert.equal(await page.evaluate(() => !!window.Clerk), false, 'a saved browser result initialized Clerk');

  await page.getByRole('link', {name: 'My Games', exact: true}).click();
  const archivePath = '/my-games/account/' + encoded + '/results';
  const resultLink = page.locator(`a.my-games-result-link[href="${archivePath}"]`);
  await resultLink.waitFor();
  await page.setViewportSize({width: 390, height: 844});
  const secondRead = untilTip(page, id);
  await resultLink.click();
  const archived = await secondRead;
  assert.equal(archived.status(), 200);
  assert.deepEqual(await archived.json(), receipt, 'room and archived result chose different tips');
  await inspectTip(page, history, receipt, 390);
  const result = page.getByRole('region', {name: 'Game result'});
  const narrow = await result.boundingBox();
  const mobileTip = await card(page).boundingBox();
  assert(mobileTip.y >= narrow.y + narrow.height - 1, 'the narrow archive should show the result then the tip');
  await page.setViewportSize({width: 1280, height: 900});
  const wide = await result.boundingBox();
  const wideTip = await card(page).boundingBox();
  assert(wideTip.x >= wide.x + wide.width - 1 && wideTip.y < wide.y + wide.height, 'the desktop archive should place the tip beside the result');
  console.log(`Saved result: ${Math.round(wideTip.x - wide.x - wide.width)}px between desktop columns; ${Math.round(mobileTip.y - narrow.y - narrow.height)}px between the stacked 390px result and tip.`);
  await capture(page, 1280);
  await page.setViewportSize({width: 320, height: 640});
  await inspectTip(page, history, receipt, 320);
  // A delayed successful tip for the old game must disappear across a rematch.
  const started = Promise.withResolvers(), release = Promise.withResolvers(), delivered = Promise.withResolvers();
  await page.route(url => pathOf(url.href) === tipPath(id), async route => {
    try {
      const response = await route.fetch();
      assert.equal(response.status(), 200);
      started.resolve();
      await release.promise;
      await route.fulfill({response});
      delivered.resolve();
    } catch (error) { started.reject(error); delivered.resolve(error); }
  }, {times: 1});
  try {
    await page.goto(roomURL);
    await started.promise;
    const rematch = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/rematch'));
    await page.getByRole('button', {name: 'Rematch', exact: true}).click();
    const response = await rematch;
    assert.equal(response.status(), 200);
    const next = await response.json();
    assert.notEqual(next.game.matchId, id);
    await page.locator('.game-table[data-turn="1"]').waitFor();
    release.resolve();
    const error = await delivered.promise;
    if (error) throw error;
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.equal(await card(page).count(), 0, 'a late tip appeared on the rematch');
    const absent = await page.request.get(tipPath(next.game.matchId), {headers: {Authorization: 'Bearer ' + identity.token}});
    assert.equal(absent.status(), 404);
    const old = await page.request.get(route, {headers: {Authorization: 'Bearer ' + identity.token}});
    assert.deepEqual(await old.json(), receipt, 'the rematch changed the original archived tip');
  } finally { release.resolve(); }
  console.log('Protected start → real finished game → My Games account results: one consistent private tip at 1280px and 390px, exact human wall and recorded draft, no guest, wrong-owner or rematch access.');
}
