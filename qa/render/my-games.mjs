// Run against the Go server and a disposable local database.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium } from 'playwright';
import { readInviteLink } from './invite-link.mjs';
import { openAllGames, openRecentGames } from './recent-games.mjs';

const base = new URL(process.env.AZUL_TEST_ORIGIN || 'http://127.0.0.1:8080');
assert(['127.0.0.1', 'localhost'].includes(base.hostname));
const evidence = process.env.AZUL_MY_GAMES_SCREENSHOTS;
const matchPath = /^\/(?:experimental\/)?room\//;
const result = page => page.getByRole('region', {name: 'Game result'});
const matches = page => page.getByRole('list', {name: 'Completed matches'}).getByRole('listitem');

async function screenshot(page, name) {
  if (!evidence) return;
  await mkdir(evidence, {recursive: true});
  await page.screenshot({path: join(evidence, `${name}.png`), fullPage: true});
}

async function openMyGames(page) {
  await page.bringToFront();
  await page.goto(base.href);
  await openAllGames(page);
}

async function readMyGames(page) {
  const response = await page.request.get('/api/my-games');
  assert.equal(response.status(), 200);
  assert.match(response.headers()['cache-control'], /no-store/);
  return (await response.json()).matches;
}

async function expectMatches(page, count) {
  await matches(page).nth(count - 1).waitFor();
  assert.equal(await matches(page).count(), count);
}

async function startTimedHuman(host, friend) {
  await host.goto(base.href);
  await host.getByRole('button', {name: /^Invite a friend/}).click();
  await host.getByRole('checkbox', {name: 'Use a chess clock'}).check();
  await host.getByLabel('Minutes per player').fill('1');
  await host.getByRole('button', {name: 'Create private game'}).click();
  await friend.goto(await readInviteLink(host));
  const started = host.waitForResponse(response => response.url().endsWith('/start') && response.request().method() === 'POST');
  await host.getByRole('button', {name: 'Start game', exact: true}).click();
  const response = await started;
  assert.equal(response.status(), 200);
  const {game} = await response.json();
  await friend.locator('.game-table').waitFor();
  return game.matchId;
}

async function roomGame(page) {
  const slug = new URL(page.url()).pathname.split('/').at(-1);
  const response = await page.request.get(`/api/rooms/${slug}`);
  assert.equal(response.status(), 200);
  const {game} = await response.json();
  assert(game, 'guest should be seated at the board');
  return game;
}

function shortRowMove(moves) {
  // Filling short pattern lines first gets a complete horizontal wall row quickly.
  return moves.reduce((best, move) =>
    move.row > 0 && (best.row === 0 || move.row < best.row) ? move : best);
}

async function finishBotGame(page) {
  let game = await roomGame(page);
  const startingRevision = game.revision;
  while (!game.finished) {
    assert.equal(game.turn, 1);
    assert(game.legalMoves.length > 0 && game.revision < startingRevision + 600,
      `bot game stalled at revision ${game.revision}`);
    const {source, color, row} = shortRowMove(game.legalMoves);
    const table = page.locator(`.game-table[data-game-revision="${game.revision}"]`);
    // Activate the actual draft controls without waiting for tile animations on each repeat.
    await table.locator(`button[data-source="${source}"][data-color="${color}"]:enabled`).first()
      .evaluate(button => button.click());
    const saved = page.waitForResponse(response => response.url().endsWith('/moves') && response.request().method() === 'POST');
    await table.locator(`.own button[data-row="${row}"]:enabled`).evaluate(button => button.click());
    const response = await saved;
    assert.equal(response.status(), 200);
    ({game} = await response.json());
  }
  await result(page).waitFor();
  return game.matchId;
}

async function playBotMatches(page, history) {
  await page.setViewportSize({width: 320, height: 568});
  await page.goto(base.href);
  await page.getByRole('button', {name: 'Beginner, computer opponent', exact: true}).click();
  assert.equal(await page.getByRole('button', {name: 'Beginner', exact: true}).getAttribute('aria-pressed'), 'true');
  const undo = page.getByRole('button', {name: 'Undo off', exact: true});
  assert.equal(await undo.getAttribute('aria-expanded'), 'false');
  await page.getByRole('button', {name: 'Master', exact: true}).scrollIntoViewIfNeeded();
  const close = page.getByRole('button', {name: 'Close computer difficulty', exact: true});
  const bounds = await close.boundingBox();
  assert(bounds && bounds.y >= 0 && bounds.y + bounds.height <= 568, 'Close stays visible while scrolling the opponent choices');
  await page.getByRole('button', {name: 'First-timer', exact: true}).click();
  await page.getByRole('button', {name: 'First-timer, computer opponent', exact: true}).waitFor();
  await page.getByRole('button', {name: 'Start game', exact: true}).click();
  await page.waitForURL(url => matchPath.test(url.pathname));
  await page.setViewportSize({width: 1280, height: 900});
  const firstRoom = page.url();
  const first = await finishBotGame(page);
  const completed = await roomGame(page);
  const scores = completed.players.map(player => player.score);
  const winner = completed.winners[0] - 1;
  assert.equal(await result(page).locator('.result-totals').innerText(), `${scores[winner]}–${scores[1 - winner]}`);
  const rematchButton = result(page).getByRole('button', {name: 'Rematch', exact: true});
  const breakdown = result(page).getByRole('table', {name: 'Scoring breakdown'});
  assert(await rematchButton.evaluate((button, table) => Boolean(button.compareDocumentPosition(table) &
    Node.DOCUMENT_POSITION_FOLLOWING), await breakdown.elementHandle()), 'Rematch precedes the score breakdown');
  await result(page).getByRole('button', {name: 'Replay match', exact: true}).click();
  const jump = page.getByRole('combobox', {name: 'Jump to', exact: true});
  for (const [label, kind] of [['Round 1 scoring', 'scoring'], ['Final scores', 'final'], ['Round 1 start', 'opening']]) {
    await jump.selectOption({label});
    await page.locator(`[data-history-kind="${kind}"]`).waitFor();
  }
  await page.getByRole('button', {name: 'Final scores', exact: true}).click();
  console.log('Completed the Classic First-timer game; checked mobile setup, score totals, rematch order and replay jumps');
  await openMyGames(history);
  assert((await readMyGames(history)).some(match => match.matchId === first));

  await result(page).getByRole('button', {name: 'Rematch', exact: true}).click();
  await page.getByRole('heading', {name: 'Round 1', exact: true}).waitFor();
  assert.equal(page.url(), firstRoom, 'solo rematch should reuse the room');
  const rematch = (await roomGame(page)).matchId;
  assert.notEqual(rematch, first);
  const active = await readMyGames(history);
  assert(active.some(match => match.matchId === first), 'rematch must preserve prior completed history');
  assert(!active.some(match => match.matchId === rematch), 'active games must stay off My Games');
  await history.bringToFront();
  await history.goto(base.href);
  const recent = await openRecentGames(history);
  const preview = `/my-games/${encodeURIComponent(first)}/replay`;
  await recent.locator(`a[href="${preview}"]`).waitFor();
  const resume = recent.locator(`a[href="${new URL(firstRoom).pathname}"]`);
  await resume.click();
  await history.waitForURL(firstRoom);
  await history.locator('.game-table').waitFor();
  assert.equal((await roomGame(history)).matchId, rematch, 'The recent-room link restores the active seat');
  assert.equal(await finishBotGame(page), rematch);
  console.log('Completed its same-room rematch');

  await page.goto(base.href);
  await page.getByRole('link', {name: 'Experimental boards'}).click();
  await page.getByRole('radio', {name: '4 × 4', exact: true}).check();
  await page.getByRole('button', {name: /Play the computer/}).click();
  await page.waitForURL(url => matchPath.test(url.pathname));
  assert.notEqual(page.url(), firstRoom, 'the new game must be in a separate room');
  const variant = await finishBotGame(page);
  assert.equal(new Set([first, rematch, variant]).size, 3);
  await page.getByRole('button', {name: 'More', exact: true}).click();
  await page.getByRole('button', {name: 'Leave game…', exact: true}).click();
  await page.getByRole('button', {name: 'Leave and close room', exact: true}).click();
  await page.waitForURL(url => url.pathname === '/experimental');
  const replay = await history.request.get(`/api/my-games/${encodeURIComponent(variant)}/replay`);
  assert.equal(replay.status(), 200, 'a completed game should remain replayable after its room closes');
  console.log('Completed the 4 × 4 Beginner game and verified its replay after closing the room');
  return {first, rematch, variant};
}

async function checkFilters(page) {
  const opponent = page.getByLabel('Opponent', {exact: true});
  await opponent.selectOption({label: 'People'});
  await expectMatches(page, 1);
  await opponent.selectOption({label: 'Bots'});
  await expectMatches(page, 3);
  const difficulty = page.getByLabel('Bot difficulty', {exact: true});
  await difficulty.selectOption({label: 'First-timer'});
  await expectMatches(page, 2);
  await difficulty.selectOption({label: 'Beginner'});
  await expectMatches(page, 1);
  await difficulty.selectOption({index: 0});
  const size = page.getByLabel('Board size', {exact: true});
  await size.selectOption({label: 'Classic (5 × 5)'});
  await expectMatches(page, 2);
  await size.selectOption({index: 0});
  await opponent.selectOption({label: 'All opponents'});
  await expectMatches(page, 4);
}

async function checkTotals(page, saved) {
  const stats = page.locator('dl[aria-label="Stats for the selected filters"]');
  const list = page.getByRole('list', {name: 'Completed matches'});
  assert.ok(await stats.evaluate((totals, games) => Boolean(games.compareDocumentPosition(totals) & Node.DOCUMENT_POSITION_FOLLOWING),
    await list.elementHandle()), 'Show replay rows before their summary stats');
  assert.deepEqual(await stats.locator('dd').allTextContents(), [
    String(saved.length),
    String(saved.filter(match => match.result === 'win').length),
    String(saved.filter(match => match.result === 'loss').length),
    String(saved.filter(match => match.result === 'tie').length),
    `${Math.round(100 * saved.filter(match => match.result === 'win').length / saved.length)}%`,
  ]);
}

async function checkReplay(owner, other, unseated, matchId) {
  const path = `/my-games/${encodeURIComponent(matchId)}/replay`;
  const replay = owner.getByRole('link', {name: 'Replay match', exact: true}).and(owner.locator(`[href="${path}"]`));
  await replay.click();
  await owner.waitForURL(url => url.pathname === path);
  await owner.getByRole('heading', {name: 'Match replay', exact: true}).waitFor();
  const ownerReplay = await owner.request.get(`/api${path}`);
  assert.equal(ownerReplay.status(), 200);
  assert.match(ownerReplay.headers()['cache-control'], /no-store/);
  const {history} = await ownerReplay.json();
  assert.equal(history.matchId, matchId);
  assert.equal(history.events[0].kind, 'opening');
  assert.equal(history.events.at(-1).kind, 'final');
  await owner.getByRole('heading', {name: 'Opening deal', exact: true}).waitFor();
  await owner.getByRole('slider', {name: 'Choose a recorded step'}).press('End');
  await owner.locator('[data-history-kind="final"]').waitFor();
  await screenshot(owner, 'my-games-replay');

  for (const visitor of [other, unseated]) {
    const response = await visitor.request.get(`/api${path}`);
    assert.equal(response.status(), 404);
    assert.match(response.headers()['cache-control'], /no-store/);
    assert(!(await response.text()).includes('"events"'));
    await visitor.goto(path);
    await visitor.getByText('This replay is unavailable in this browser.', {exact: true}).waitFor();
    assert.equal(await visitor.getByRole('slider').count(), 0);
    assert.equal(await visitor.locator('[data-live-coach], [data-explain-move]').count(), 0);
  }
}

const browser = await chromium.launch({executablePath: process.env.CHROMIUM_EXECUTABLE});
try {
  const owner = await browser.newContext({viewport: {width: 1280, height: 900}, baseURL: base.href, locale: 'en-US'});
  const friend = await browser.newContext({baseURL: base.href});
  const unseated = await browser.newContext({baseURL: base.href});
  const [history, play, human, opponent, outsider] = await Promise.all([
    owner.newPage(), owner.newPage(), owner.newPage(), friend.newPage(), unseated.newPage(),
  ]);
  for (const page of [history, play, human, opponent, outsider]) page.setDefaultTimeout(15000);
  await history.bringToFront();
  await history.goto(base.href);
  const writes = [];
  const observe = request => { if (request.method() !== 'GET') writes.push(request.method()); };
  history.on('request', observe);
  const recent = await openRecentGames(history);
  await recent.getByText('No recent games yet.', {exact: true}).waitFor();
  assert.deepEqual(writes, [], 'Fresh browser menu must not create a guest or a game');
  assert.deepEqual(await owner.cookies(), [], 'Opening an empty menu must not issue a browser credential');
  history.off('request', observe);
  await openMyGames(history);
  await history.getByText('No completed games yet.', {exact: true}).waitFor();
  assert.deepEqual(await readMyGames(history), []);
  const humanMatch = await startTimedHuman(human, opponent);
  const {first, rematch, variant} = await playBotMatches(play, history);
  await Promise.all([human, opponent].map(page => result(page).waitFor({timeout: 75000})));
  const friendGames = await readMyGames(opponent);
  assert.equal(friendGames.length, 1);
  assert.equal(friendGames[0].matchId, humanMatch);

  await openMyGames(history);
  const saved = await readMyGames(history);
  assert.deepEqual(new Set(saved.map(match => match.matchId)), new Set([first, rematch, variant, humanMatch]));
  assert.equal(saved.length, 4, 'each completed match should appear once');
  assert(saved.every(match => match.replayAvailable));
  assert.deepEqual([saved.find(match => match.matchId === humanMatch).result, friendGames[0].result].sort(), ['loss', 'win']);
  assert.deepEqual(saved.filter(match => match.opponentType === 'bot').map(match => match.boardSize).sort(), [4, 5, 5]);
  await expectMatches(history, 4);
  await checkTotals(history, saved);
  await screenshot(history, 'my-games-desktop');
  await checkFilters(history);
  await history.goto(base.href);
  const completed = await openRecentGames(history);
  const replayRows = completed.locator('a[href^="/my-games/"]');
  await replayRows.nth(2).waitFor();
  assert.deepEqual(await replayRows.evaluateAll(links => links.map(link => link.getAttribute('href'))),
    saved.slice(0, 3).map(match => `/my-games/${encodeURIComponent(match.matchId)}/replay`),
    'Recent games shows the newest three completed matches');
  await history.goto('/my-games');
  await history.reload();
  await expectMatches(history, 4);
  assert.deepEqual(await readMyGames(history), saved);
  console.log('Four completions survived rematch and reload across three rooms; all three filters returned matching games');

  const cookies = await owner.cookies();
  const roomCookie = cookies.find(cookie => cookie.name === 'azul_guest_local');
  const historyCookie = cookies.find(cookie => cookie.name === 'azul_history_local');
  assert(roomCookie?.httpOnly && historyCookie?.httpOnly);
  assert.equal(historyCookie.sameSite, 'Lax');
  assert(historyCookie.expires > roomCookie.expires);
  await owner.clearCookies({name: 'azul_guest_local'});
  await history.reload();
  await expectMatches(history, 4);
  assert.deepEqual(await readMyGames(history), saved, 'history cookie must survive removal of room-seat cookie');

  await history.setViewportSize({width: 320, height: 700});
  assert(await history.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
    'My Games should fit a 320px viewport');
  await screenshot(history, 'my-games-mobile');
  await checkReplay(history, opponent, outsider, first);
  await openMyGames(outsider);
  await outsider.getByText('No completed games yet.', {exact: true}).waitFor();
  assert.deepEqual(await readMyGames(outsider), []);
  console.log('A seat-cookie reset retained My Games; another guest and an unseated context could not read a private replay');
} finally {
  await browser.close();
}
