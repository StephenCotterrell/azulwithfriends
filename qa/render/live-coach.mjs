// Run against the built frontend and a disposable local Go server/database.
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium } from 'playwright';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname), 'use a disposable local server');
const practice = page => page.getByRole('button', {name: 'Practice with coach', exact: true});
const report = page => page.locator('[data-live-coach-report]');
const botResult = page => page.locator('[data-live-bot-result]');
const sameMove = (a, b) => a.source === b.source && a.color === b.color && a.row === b.row;

async function json(response, expected = 200) {
  if (response.status() !== expected) assert.fail(`${response.url()}: HTTP ${response.status()} ${await response.text()}`);
  return response.json();
}

async function setup(page, level) {
  await page.goto(base.href);
  await page.locator('.entry-solo').click();
  await page.locator(`label:has(input[value="${level}"])`).click();
  await page.getByLabel('Undo', {exact: true}).selectOption('unlimited');
  const created = page.waitForResponse(r => r.url().endsWith('/api/solo-games') && r.request().method() === 'POST');
  await page.getByRole('button', {name: /^Start against /}).click();
  assert.equal((await created).status(), 201);
  await page.waitForURL(url => url.origin === base.origin && url.pathname.startsWith('/room/'));
  await practice(page).waitFor();
  assert.equal(await report(page).count(), 0, 'a fresh game disclosed the pick before the user opted in');
  return new URL(`/api/rooms/${new URL(page.url()).pathname.split('/').at(-1)}`, base).href;
}

async function snapshot(page, path) {
  const [room, history] = await Promise.all([path, `${path}/history`].map(async url => json(await page.request.get(url))));
  return {room, history};
}

async function selectPrediction(page, move) {
  await page.locator('[data-coach-prediction-source]').selectOption(`${move.source}:${move.color}`);
  const rows = page.locator('[data-coach-prediction-row]');
  assert.equal(await rows.inputValue(), '', 'a tile group preselected a destination');
  await rows.selectOption(String(move.row));
}

async function revealConfiguredBot(page, game, level) {
  const response = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/bot-pick') && r.request().method() === 'POST');
  await page.getByRole('button', {name: 'What would this bot play?', exact: true}).click();
  const returned = await response;
  assert.deepEqual(returned.request().postDataJSON(), {matchId: game.matchId, revision: game.revision});
  const bot = await json(returned);
  assert.equal(bot.difficulty, level);
  assert.equal(bot.matchId, game.matchId);
  assert.equal(bot.revision, game.revision);
  assert(game.legalMoves.some(move => sameMove(move, bot.move)));
  await botResult(page).waitFor();
  const text = (await botResult(page).innerText()).toLowerCase();
  assert(text.includes(level), text);
  const {source, color, row} = bot.move;
  const supply = source ? game.factories[source - 1] : game.center;
  const count = supply.filter(tile => tile === color).length;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  assert(text.includes(`would take ${count} ${color} from ${from} → ${to}`), text);
  return bot.move;
}

async function checkAgreement(page, coach, bot) {
  const expected = sameMove(coach, bot) ? 'matches' : 'differs from';
  const agreement = page.locator('[data-live-coach-agreement]');
  await agreement.waitFor();
  assert.equal(await agreement.innerText(), `This move ${expected} the coach’s pick.`);
  return expected;
}

async function reveal(page, game, prediction) {
  const response = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/coach') && r.request().method() === 'POST');
  await page.locator('[data-coach-reveal]').click();
  const received = await response;
  assert.deepEqual(received.request().postDataJSON(), {matchId: game.matchId, revision: game.revision, ...(prediction && {prediction})});
  const data = await json(received);
  assert.equal(data.matchId, game.matchId);
  assert.equal(data.revision, game.revision);
  assert.equal(data.round, game.round);
  await report(page).waitFor();
  const pickCard = report(page).locator('[data-coach-branch="pick"]');
  await pickCard.getByRole('heading', {name: 'Coach’s pick', exact: true}).waitFor();
  await checkBranch(pickCard, data.pick);
  await checkReply(pickCard, data.replyToPick);
  const predicted = report(page).locator('[data-coach-branch="prediction"]');
  if (prediction && !sameMove(prediction, data.pick.move)) {
    assert.deepEqual(data.prediction.move, prediction);
    await predicted.getByRole('heading', {name: 'Your prediction', exact: true}).waitFor();
    await checkBranch(predicted, data.prediction);
    await checkReply(predicted, data.replyToPrediction);
  } else {
    assert.equal(await predicted.count(), 0, 'empty or matching guess was rendered as another move');
    if (prediction) assert.match(await report(page).innerText(), /prediction matches/i);
  }
  const alternatives = report(page).locator('[data-coach-branch="alternative"]');
  assert.equal(await alternatives.count(), data.alternatives.length);
  for (const [i, alt] of data.alternatives.entries()) {
    const card = alternatives.nth(i);
    await card.getByRole('heading', {name: `Alternative ${i + 1}`, exact: true}).waitFor();
    await checkBranch(card, alt);
  }
  return data;
}

async function checkBranch(card, branch) {
  const text = (await card.innerText()).replace(/\s+/g, ' ');
  const {source, color, row} = branch.move;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  assert(text.includes(`${branch.taken} ${color} from ${from} → ${to}`), text);
  const points = branch.roundEnded ? branch.awarded : branch.ifScoredNow;
  assert(text.includes(`+${points.wall} wall · ${points.penalty ? `−${points.penalty} floor` : 'no floor penalty'}`), text);
  assert(text.includes(branch.roundEnded ? `If played · ${branch.gameEnded ? 'Final' : 'Round-end'} score ${branch.scoreAfter} from ${branch.scoreBefore}` : 'If played and scored now'), text);
}

async function checkReply(card, reply) {
  const label = card.getByText('Possible bot reply', {exact: true});
  if (!reply) return assert.equal(await label.count(), 0);
  await label.waitFor();
  const {source, row, color} = reply.move;
  const from = source ? `factory ${source}` : 'center';
  const to = row ? `line ${row}` : 'floor';
  const text = (await card.innerText()).replace(/\s+/g, ' ');
  assert(text.includes(`Possible bot reply · ${reply.taken} ${color} from ${from} → ${to}`), text);
}

async function freshOpen(page) {
  await page.reload();
  await practice(page).click();
  assert.equal(await page.locator('[data-coach-prediction-source]').inputValue(), '');
  assert.equal(await report(page).count(), 0, 'opening practice should not disclose the pick');
}

async function capture(page, width) {
  const card = report(page);
  const bounds = await card.evaluate(element => {
    const {left, right} = element.getBoundingClientRect();
    return {left, right, docWidth: document.documentElement.scrollWidth, overflow: element.scrollWidth - element.clientWidth};
  });
  assert.equal(bounds.docWidth, width, 'expanded coach widened the mobile page');
  assert(bounds.left >= -1 && bounds.right <= width + 1 && bounds.overflow <= 1, JSON.stringify(bounds));
  if (process.env.AZUL_COACH_SCREENSHOTS) {
    await mkdir(process.env.AZUL_COACH_SCREENSHOTS, {recursive: true});
    await card.evaluate(element => element.scrollIntoView({block: 'start'}));
    await page.screenshot({path: join(process.env.AZUL_COACH_SCREENSHOTS, `live-coach-${width}.png`)});
    await botResult(page).evaluate(element => element.scrollIntoView({block: 'center'}));
    await page.screenshot({path: join(process.env.AZUL_COACH_SCREENSHOTS, `live-opponent-${width}.png`)});
  }
}

async function undoDuringReveal(page, game) {
  const received = Promise.withResolvers();
  const release = Promise.withResolvers();
  const delivered = Promise.withResolvers();
  await page.route('**/api/rooms/*/coach', async route => {
    try {
      const response = await route.fetch();
      const advice = await json(response);
      assert.equal(advice.revision, game.revision);
      received.resolve();
      await release.promise;
      await route.fulfill({response});
    } catch (error) {
      received.reject(error);
      throw error;
    } finally { delivered.resolve(); }
  }, {times: 1});
  try {
    await page.locator('[data-coach-reveal]').click();
    await received.promise;
    const undone = page.waitForResponse(r => r.url().endsWith('/undo') && r.request().method() === 'POST');
    await page.getByRole('button', {name: 'Undo', exact: true}).click();
    const restored = await json(await undone);
    await page.locator(`[data-game-revision="${restored.game.revision}"]`).waitFor();
    release.resolve();
    await delivered.promise;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    return restored.game;
  } finally { release.resolve(); }
}

async function testSolo(browser, width, height) {
  const page = await browser.newPage({viewport: {width, height}, isMobile: true, hasTouch: true});
  page.setDefaultTimeout(8000);
  try {
    let calls = 0, botCalls = 0, moves = 0;
    page.on('request', request => {
      const path = new URL(request.url()).pathname;
      if (path.endsWith('/coach')) calls++;
      if (path.endsWith('/bot-pick')) botCalls++;
      if (path.endsWith('/moves')) moves++;
    });
    const level = width === 320 ? 'beginner' : 'competitive';
    const path = await setup(page, level);
    const initial = await snapshot(page, path);
    const game = initial.room.game;
    await practice(page).click();
    assert.equal(await report(page).count(), 0);
    assert.equal(calls, 0, 'starting a match or opening practice requested a hint implicitly');
    assert.equal(botCalls, 0, 'the opponent was queried without an explicit reveal');
    const bot = await revealConfiguredBot(page, game, level);
    assert.equal(calls, 0, 'asking about the configured opponent revealed the coach');
    assert.equal(moves, 0, 'the opponent reveal submitted a draft');
    assert.equal(await report(page).count(), 0);
    assert.equal(await page.locator('[data-live-coach-agreement]').count(), 0);
    assert.deepEqual(await snapshot(page, path), initial, 'the opponent reveal changed the room or history');
    const direct = await reveal(page, game);
    assert.equal(calls, 1);
    assert.equal(botCalls, 1, 'revealing the coach also requested the opponent');
    const agreement = await checkAgreement(page, direct.pick.move, bot);
    if (level === 'competitive') assert(sameMove(direct.pick.move, bot), 'Competitive and the coach should pick the same deterministic move');
    assert(game.legalMoves.some(move => sameMove(move, direct.pick.move)), 'revealed pick is not legal');
    assert.equal(direct.prediction, undefined);
    assert.deepEqual(await snapshot(page, path), initial, 'direct reveal changed the game or recorded history');

    await freshOpen(page);
    // Keep a different tile group selected on the real board while choosing a
    // full independent guess inside the coach. A normal placement should still work.
    const guess = game.legalMoves.find(move => move.row === 0 && !sameMove(move, direct.pick.move));
    const played = game.legalMoves.find(move => move.row > 0 && (move.source !== guess.source || move.color !== guess.color));
    assert(guess && played);
    const realTile = page.locator(`.tile-group[data-source="${played.source}"][data-color="${played.color}"]`).first();
    await realTile.click();
    await selectPrediction(page, guess);
    assert.equal(calls, 1, 'choosing a prediction revealed the coach pick');
    const compared = await reveal(page, game, guess);
    assert.deepEqual(compared.pick.move, direct.pick.move);
    assert.equal(botCalls, 1, 'submitting a prediction also requested the opponent');
    assert.equal(await botResult(page).count(), 0, 'reopening practice retained a prior opponent answer');
    const secondBot = await revealConfiguredBot(page, game, level);
    assert.deepEqual(secondBot, bot);
    await checkAgreement(page, compared.pick.move, secondBot);
    assert.equal(moves, 0);
    assert.equal(await realTile.getAttribute('aria-pressed'), 'true', 'practice overwrote a real board selection');
    assert.deepEqual(await snapshot(page, path), initial, 'comparing a prediction changed the room or history');
    await capture(page, width);

    const saved = page.waitForResponse(r => r.url().endsWith('/moves') && r.request().method() === 'POST');
    await page.locator(`.own button[data-row="${played.row}"]`).click();
    const after = await json(await saved);
    await page.locator(`[data-game-revision="${after.game.revision}"]`).waitFor();
    assert(after.game.revision > game.revision);
    assert.equal(await report(page).count(), 0, 'old report survived playing a draft');
    assert.equal(await botResult(page).count(), 0, 'opponent pick survived playing a draft');
    await practice(page).click();
    await revealConfiguredBot(page, after.game, level);
    const restored = await undoDuringReveal(page, after.game);
    assert(restored.revision > after.game.revision);
    assert.equal(await report(page).count(), 0, 'old report survived undo');
    assert.equal(await botResult(page).count(), 0, 'old opponent pick survived undo');
    await practice(page).click();
    await selectPrediction(page, direct.pick.move);
    await reveal(page, restored, direct.pick.move);
    console.log(`${width}px: ${level} ${agreement} the coach. Independent reveals, predictions, normal move and undo verified against the local API`);

    if (width === 320) {
      // The server commits automatic bot drafts before returning control. Hold
      // a bot-turn public frame in this browser to check its transitional UI.
      await page.route('**/api/rooms/*', async route => {
        const response = await route.fetch();
        const room = await response.json();
        room.game.turn = 2;
        room.game.legalMoves = [];
        await route.fulfill({response, json: room});
      });
      await page.reload();
      await page.locator('.game-table[data-turn="2"]').waitFor();
      assert.equal(await page.locator('[data-live-coach]').count(), 0, 'bot turn exposed human practice');
    }
  } finally { await page.close(); }
}

async function testUnsupportedGames(browser) {
  const host = await browser.newPage();
  const guest = await browser.newPage();
  try {
    await host.goto(base.href);
    await host.locator('.entry-create').click();
    await host.getByRole('button', {name: 'Create private game'}).click();
    await guest.goto(await host.locator('#invite-link').inputValue());
    await host.getByRole('button', {name: 'Start game', exact: true}).click();
    for (const page of [host, guest]) {
      await page.locator('.game-table').waitFor();
      assert.equal(await page.locator('[data-live-coach]').count(), 0);
    }
    console.log('Both seats of a real two-player game had no live coach');
    const variant = await json(await host.request.post(new URL('/api/solo-games', base).href, {
      data: {id: randomUUID(), level: 'beginner', variant: 4},
    }), 201);
    await host.goto(new URL(`/experimental/room/${variant.slug}`, base).href);
    await host.locator('.game-table[data-variant="4"][data-turn="1"]').waitFor();
    assert.equal(await host.locator('[data-live-coach]').count(), 0, 'the experimental board exposed Classic coaching');
    console.log('The real four-color game kept its normal drafting controls without a coach');
  } finally { await Promise.all([host.close(), guest.close()]); }
}

const browser = await chromium.launch({executablePath: process.env.CHROMIUM_EXECUTABLE});
try {
  await testSolo(browser, 320, 640);
  await testSolo(browser, 375, 812);
  await testUnsupportedGames(browser);
} finally { await browser.close(); }
